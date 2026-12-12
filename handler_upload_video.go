package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/database"
	"github.com/google/uuid"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

func (cfg *apiConfig) handlerUploadVideo(w http.ResponseWriter, r *http.Request) {
	//prendo il file (come io.ReadCloser) dalla request con un massimo di 1GB
	r.Body = http.MaxBytesReader(w, r.Body, 1<<30)

	//Ottengo il video ID (sia stiìringato che come uuid) dal URL
	videoIDString := r.PathValue("videoID")
	videoID, err := uuid.Parse(videoIDString)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid video ID: ", err)
		return
	}

	//autentico lo user
	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't find JWT", err)
		return
	}

	userID, err := auth.ValidateJWT(token, cfg.jwtSecret)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't validate JWT", err)
		return
	}

	fmt.Println("uploading video for ", videoID, "by user", userID)

	//prendo i meta dati del video dal database
	//e returno un errore se lo user della richiesta non è il proprietario del video
	videoDB, err := cfg.db.GetVideo(videoID)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Video doesn't exists", err)
		return
	}
	if videoDB.UserID != userID {
		respondWithError(w, http.StatusUnauthorized, "Video doesn't exists", err)
		return
	}

	//metto in RAM i file e gli header
	file, header, err := r.FormFile("video")
	if err != nil {
		respondWithError(w, 500, "Failed to extract the video file", err)
		return
	}
	defer file.Close()

	//estarggo i mediaType e verifico che siano mp4
	mediaType, _, err := mime.ParseMediaType(header.Header.Get("Content-Type"))
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid media type", err)
		return
	}
	if mediaType != "video/mp4" {
		respondWithError(w, http.StatusBadRequest, "Invalid media type", err)
		return
	}

	//salvo temporaneamente il file su disco
	fileDisco, err := os.CreateTemp("", "tubely-upload.mp4")
	if err != nil {
		respondWithError(w, 500, "Error during the creation of the file in the disk: ", err)
		return
	}
	defer os.Remove(fileDisco.Name())
	defer fileDisco.Close()
	_, err = io.Copy(fileDisco, file)
	if err != nil {
		respondWithError(w, 500, "Error copying the file on disk: ", err)
		return
	}
	fileDisco.Seek(0, io.SeekStart)

	//calcolo l'aspect ratio
	aspectRatio, err := getVideoAspectRatio(fileDisco.Name())
	if err != nil {
		respondWithError(w, 500, "Error getting the aspect ratio of the video: ", err)
		return
	}
	switch aspectRatio {
	case "16:9":
		aspectRatio = "landscape"
	case "9:16":
		aspectRatio = "portrait"
	}

	//creo il file con il moove atom all'inizio per il faststart
	filepath, err := processVideoForFastStart(fileDisco.Name())
	if err != nil {
		respondWithError(w, 500, "Error creating the temporary faststart file: ", err)
		return
	}
	fileDiscoFastStart, err := os.Open(filepath)
	if err != nil {
		respondWithError(w, 500, "Error opening the faststart file: ", err)
		return
	}
	defer os.Remove(fileDiscoFastStart.Name())
	defer fileDiscoFastStart.Close()

	//carico il file nel bucket dell's3
	bucketName := cfg.s3Bucket

	numero_casuale := make([]byte, 32)
	rand.Read(numero_casuale)
	nome_file := aspectRatio + "/" + base64.RawURLEncoding.EncodeToString(numero_casuale) + ".mp4"

	input := s3.PutObjectInput{
		Bucket:      &bucketName,
		Key:         &nome_file,
		Body:        fileDiscoFastStart,
		ContentType: &mediaType,
	}

	_, err = cfg.s3Client.PutObject(context.Background(), &input)
	if err != nil {
		respondWithError(w, 500, "Error putting the file in s3: ", err)
		return
	}

	//modifico il videoURL nel database, attraverso un signed URL per accedere agli oggetti del bucket privato
	url := fmt.Sprintf("%s,%s", cfg.s3Bucket, nome_file)
	videoDB.VideoURL = &url
	err = cfg.db.UpdateVideo(videoDB)
	if err != nil {
		respondWithError(w, 500, "Error updating the video URL in database: ", err)
		return
	}
}

func getVideoAspectRatio(filepath string) (string, error) {
	//structs per i json
	type streams struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	type aspectRatio struct {
		Streams []streams `json:"streams"`
	}

	//eseguo il comando
	comando := exec.Command("ffprobe", "-v", "error", "-print_format", "json", "-show_streams", filepath) //creao il comando
	buffer := bytes.Buffer{}                                                                              //creao il buffer in cui inserire l'output
	comando.Stdout = &buffer                                                                              //scirvo dove inserire l'output
	err := comando.Run()                                                                                  //runno il comando
	if err != nil {
		return "", fmt.Errorf("error running comand")
	}

	//codifico il json nella struct ed ottengo la lunghezza e la larghezza
	asRatio := aspectRatio{}
	err = json.Unmarshal(buffer.Bytes(), &asRatio)
	if err != nil {
		return "", err
	}

	if len(asRatio.Streams) == 0 {
		return "", fmt.Errorf("no streams found")
	}
	lunghezza := asRatio.Streams[0].Width
	altezza := asRatio.Streams[0].Height

	//calcolo il ratio
	ratioStr := ""
	ratio := float64(lunghezza) / float64(altezza)
	if ratio > 1.7 && ratio < 1.8 {
		ratioStr = "16:9"
	} else if ratio > 0.5 && ratio < 0.6 {
		ratioStr = "9:16"
	} else {
		ratioStr = "other"
	}

	return ratioStr, nil
}

func processVideoForFastStart(filepath string) (string, error) {
	new_filepath := filepath + ".processing"

	command := exec.Command("ffmpeg", "-i", filepath, "-c", "copy", "-movflags", "faststart", "-f", "mp4", new_filepath)
	err := command.Run()
	if err != nil {
		return "", err
	}

	return new_filepath, nil
}

func generatePresignedURL(s3Client *s3.Client, bucket, key string, expireTime time.Duration) (string, error) {
	presignClient := s3.NewPresignClient(s3Client)
	input := s3.GetObjectInput{
		Bucket: &bucket,
		Key:    &key,
	}
	oggetto, err := presignClient.PresignGetObject(context.Background(), &input, s3.WithPresignExpires(expireTime))
	if err != nil {
		return "", err
	}

	return oggetto.URL, nil
}

func (cfg *apiConfig) dbVideoToSignedVideo(video database.Video) (database.Video, error) {
	if video.VideoURL == nil {
		return video, nil
	}
	videoURL := *(video.VideoURL)
	metaDati := strings.Split(videoURL, ",")
	if len(metaDati) != 2 {
		return video, fmt.Errorf("Error in the bucket,key URL")
	}
	bucket := metaDati[0]
	key := metaDati[1]

	videoURL, err := generatePresignedURL(cfg.s3Client, bucket, key, time.Minute*5)
	if err != nil {
		return video, err
	}

	video.VideoURL = &videoURL
	return video, nil
}
